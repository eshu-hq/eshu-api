// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package suppression

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/factmeta"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	lockstore "github.com/eshu-hq/eshu-api/internal/pgstore/lock"
	"github.com/eshu-hq/eshu-api/internal/pgstore/wake"
)

type recordedSQLCall struct {
	method string
	query  string
	args   []any
}

type stubSQLResult struct {
	rowsAffected int64
	err          error
}

func (r stubSQLResult) LastInsertId() (int64, error) { return 0, nil }
func (r stubSQLResult) RowsAffected() (int64, error) { return r.rowsAffected, r.err }

type stubRows struct {
	values [][]any
	idx    int
	err    error
}

func (r *stubRows) Next() bool {
	if r.idx >= len(r.values) {
		return false
	}
	r.idx++
	return true
}

func (r *stubRows) Scan(dest ...any) error {
	row := r.values[r.idx-1]
	for i := range dest {
		switch ptr := dest[i].(type) {
		case *string:
			*ptr = row[i].(string)
		}
	}
	return nil
}

func (r *stubRows) Err() error   { return r.err }
func (r *stubRows) Close() error { return nil }

type recordingExecQueryer struct {
	calls       []recordedSQLCall
	execResults []sql.Result
	execErrs    []error
	queryRows   []db.Rows
	queryErrs   []error
}

func (r *recordingExecQueryer) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	idx := 0
	for _, c := range r.calls {
		if c.method == "exec" {
			idx++
		}
	}
	r.calls = append(r.calls, recordedSQLCall{method: "exec", query: query, args: args})
	if idx < len(r.execErrs) && r.execErrs[idx] != nil {
		return nil, r.execErrs[idx]
	}
	if idx < len(r.execResults) && r.execResults[idx] != nil {
		return r.execResults[idx], nil
	}
	return stubSQLResult{rowsAffected: 1}, nil
}

func (r *recordingExecQueryer) QueryContext(_ context.Context, query string, args ...any) (db.Rows, error) {
	idx := 0
	for _, c := range r.calls {
		if c.method == "query" {
			idx++
		}
	}
	r.calls = append(r.calls, recordedSQLCall{method: "query", query: query, args: args})
	if idx < len(r.queryErrs) && r.queryErrs[idx] != nil {
		return nil, r.queryErrs[idx]
	}
	if idx < len(r.queryRows) && r.queryRows[idx] != nil {
		return r.queryRows[idx], nil
	}
	return &stubRows{}, nil
}

func TestUpsertStreamingFactsIncludesIngestedAtAndUpstreamConflictGuard(t *testing.T) {
	t.Parallel()

	loc := time.FixedZone("EST", -5*3600)
	observedLocal := time.Date(2026, 4, 15, 10, 30, 0, 123456000, loc)
	wantUTC := observedLocal.UTC()

	rec := &recordingExecQueryer{
		queryRows: []db.Rows{&stubRows{values: [][]any{{"suppression_fact_abc"}}}},
	}
	stream := make(chan factmeta.Envelope, 1)
	stream <- factmeta.Envelope{
		FactID:           "suppression_fact_abc",
		ScopeID:          vulnerabilitySuppressionScopeID,
		GenerationID:     "suppression_gen_1",
		FactKind:         factmeta.VulnerabilitySuppressionFactKind,
		StableFactKey:    "supp-1",
		SchemaVersion:    factmeta.VulnerabilitySuppressionSchemaVersionV1,
		CollectorKind:    "vulnerability_intelligence",
		FencingToken:     42,
		SourceConfidence: factmeta.SourceConfidenceReported,
		ObservedAt:       observedLocal,
		IsTombstone:      false,
		Payload:          map[string]any{"suppression_id": "supp-1"},
		SourceRef: factmeta.Ref{
			SourceSystem: "eshu_policy",
			ScopeID:      vulnerabilitySuppressionScopeID,
			GenerationID: "suppression_gen_1",
			FactKey:      "supp-1",
		},
	}
	close(stream)

	stats, err := upsertStreamingFacts(
		context.Background(),
		rec,
		stream,
		vulnerabilitySuppressionScopeID,
		"suppression_gen_1",
		nil,
	)
	if err != nil {
		t.Fatalf("upsertStreamingFacts error: %v", err)
	}
	if stats.Rows != 1 || stats.Batches != 1 {
		t.Fatalf("stats = %+v, want {Rows:1 Batches:1}", stats)
	}
	if len(rec.calls) != 1 {
		t.Fatalf("got %d SQL calls, want 1", len(rec.calls))
	}

	call := rec.calls[0]
	for _, wantFrag := range []string{
		"INSERT INTO fact_records",
		"observed_at, ingested_at, is_tombstone, payload, domain_family",
		"$17::jsonb, $18",
		"ON CONFLICT (domain_family, fact_id) DO UPDATE SET",
		"ingested_at = EXCLUDED.ingested_at",
		"observed_at = EXCLUDED.observed_at",
		"WHERE fact_records.fencing_token <= EXCLUDED.fencing_token",
		"AND fact_records.scope_id = EXCLUDED.scope_id",
		"AND fact_records.generation_id = EXCLUDED.generation_id",
		"fact_records.payload IS DISTINCT FROM EXCLUDED.payload",
		"RETURNING fact_id",
	} {
		if !strings.Contains(call.query, wantFrag) {
			t.Errorf("upsert SQL missing %q;\ngot:\n%s", wantFrag, call.query)
		}
	}

	if len(call.args) != 18 {
		t.Fatalf("got %d bound parameters, want 18", len(call.args))
	}
	if got := call.args[0]; got != "suppression_fact_abc" {
		t.Errorf("arg[0] (fact_id) = %v, want suppression_fact_abc", got)
	}
	if got := call.args[1]; got != vulnerabilitySuppressionScopeID {
		t.Errorf("arg[1] (scope_id) = %v, want %s", got, vulnerabilitySuppressionScopeID)
	}
	if got := call.args[2]; got != "suppression_gen_1" {
		t.Errorf("arg[2] (generation_id) = %v, want suppression_gen_1", got)
	}
	if got := call.args[3]; got != factmeta.VulnerabilitySuppressionFactKind {
		t.Errorf("arg[3] (fact_kind) = %v, want %s", got, factmeta.VulnerabilitySuppressionFactKind)
	}
	if got := call.args[4]; got != "supp-1" {
		t.Errorf("arg[4] (stable_fact_key) = %v, want supp-1", got)
	}
	if got := call.args[5]; got != factmeta.VulnerabilitySuppressionSchemaVersionV1 {
		t.Errorf("arg[5] (schema_version) = %v, want %s", got, factmeta.VulnerabilitySuppressionSchemaVersionV1)
	}
	if got := call.args[6]; got != "vulnerability_intelligence" {
		t.Errorf("arg[6] (collector_kind) = %v, want vulnerability_intelligence", got)
	}
	if got := call.args[7]; got != int64(42) {
		t.Errorf("arg[7] (fencing_token) = %v, want 42", got)
	}
	if got := call.args[8]; got != factmeta.SourceConfidenceReported {
		t.Errorf("arg[8] (source_confidence) = %v, want %s", got, factmeta.SourceConfidenceReported)
	}
	if got := call.args[9]; got != "eshu_policy" {
		t.Errorf("arg[9] (source_system) = %v, want eshu_policy", got)
	}
	if got := call.args[10]; got != "supp-1" {
		t.Errorf("arg[10] (source_fact_key) = %v, want supp-1", got)
	}
	if got := call.args[11]; got != nil {
		t.Errorf("arg[11] (source_uri) = %#v, want nil", got)
	}
	if got := call.args[12]; got != nil {
		t.Errorf("arg[12] (source_record_id) = %#v, want nil", got)
	}
	gotObserved, ok := call.args[13].(time.Time)
	if !ok || !gotObserved.Equal(wantUTC) || gotObserved.Location() != time.UTC {
		t.Errorf("arg[13] (observed_at) = %v (%v), want %v UTC", call.args[13], gotObserved.Location(), wantUTC)
	}
	gotIngested, ok := call.args[14].(time.Time)
	if !ok || !gotIngested.Equal(wantUTC) || gotIngested.Location() != time.UTC {
		t.Errorf("arg[14] (ingested_at) = %v (%v), want %v UTC", call.args[14], gotIngested.Location(), wantUTC)
	}
	if got := call.args[15]; got != false {
		t.Errorf("arg[15] (is_tombstone) = %v, want false", got)
	}
	payloadBytes, ok := call.args[16].([]byte)
	if !ok || string(payloadBytes) != `{"suppression_id":"supp-1"}` {
		t.Errorf("arg[16] (payload) = %#v, want json bytes", call.args[16])
	}
	if got := call.args[17]; got != string(factmeta.DomainFamilySupplyChain) {
		t.Errorf("arg[17] (domain_family) = %v, want %s", got, factmeta.DomainFamilySupplyChain)
	}
}

func TestUpsertStreamingFactsValidationAndDefaults(t *testing.T) {
	t.Parallel()

	if _, err := upsertStreamingFacts(context.Background(), nil, nil, "s", "g", nil); err == nil {
		t.Fatal("nil database: got nil error, want error")
	}
	stats, err := upsertStreamingFacts(context.Background(), &recordingExecQueryer{}, nil, "s", "g", nil)
	if err != nil || stats.Rows != 0 || stats.Batches != 0 {
		t.Fatalf("nil stream: got (%+v, %v), want zero stats and nil error", stats, err)
	}

	now := time.Date(2026, 4, 15, 15, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		env  factmeta.Envelope
	}{
		{
			name: "scope mismatch",
			env: factmeta.Envelope{
				FactID: "f1", ScopeID: "other", GenerationID: "g1",
				FactKind: factmeta.VulnerabilitySuppressionFactKind, ObservedAt: now,
			},
		},
		{
			name: "generation mismatch",
			env: factmeta.Envelope{
				FactID: "f1", ScopeID: "s1", GenerationID: "other",
				FactKind: factmeta.VulnerabilitySuppressionFactKind, ObservedAt: now,
			},
		},
		{
			name: "zero observed_at",
			env: factmeta.Envelope{
				FactID: "f1", ScopeID: "s1", GenerationID: "g1",
				FactKind: factmeta.VulnerabilitySuppressionFactKind,
			},
		},
		{
			name: "invalid source_confidence",
			env: factmeta.Envelope{
				FactID: "f1", ScopeID: "s1", GenerationID: "g1",
				FactKind: factmeta.VulnerabilitySuppressionFactKind, ObservedAt: now,
				SourceConfidence: "bogus",
			},
		},
		{
			name: "unknown fact_kind",
			env: factmeta.Envelope{
				FactID: "f1", ScopeID: "s1", GenerationID: "g1",
				FactKind: "not.a.real.kind", ObservedAt: now,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ch := make(chan factmeta.Envelope, 1)
			ch <- tc.env
			close(ch)
			if _, err := upsertStreamingFacts(context.Background(), &recordingExecQueryer{}, ch, "s1", "g1", nil); err == nil {
				t.Fatalf("%s: expected error, got nil", tc.name)
			}
		})
	}

	// Verify defaults match upstream guardedFactValuesFor when optional fields are empty.
	rec := &recordingExecQueryer{}
	ch := make(chan factmeta.Envelope, 1)
	ch <- factmeta.Envelope{
		FactID:       "f-default",
		ScopeID:      "s1",
		GenerationID: "g1",
		FactKind:     factmeta.VulnerabilitySuppressionFactKind,
		ObservedAt:   now,
		SourceRef:    factmeta.Ref{SourceSystem: "eshu_policy", FactKey: "k1"},
	}
	close(ch)
	if _, err := upsertStreamingFacts(context.Background(), rec, ch, "s1", "g1", nil); err != nil {
		t.Fatalf("defaulted envelope error: %v", err)
	}
	args := rec.calls[0].args
	if args[5] != "0.0.0" || args[6] != "eshu_policy" || args[8] != "unknown" {
		t.Fatalf("defaults = (schema=%v collector=%v confidence=%v), want (0.0.0, eshu_policy, unknown)", args[5], args[6], args[8])
	}
}

func TestUpsertStreamingFactsZeroReturnedRowsDoesNotAdvanceStats(t *testing.T) {
	t.Parallel()

	// Empty stubRows simulates an ON CONFLICT DO UPDATE filtered out by the
	// fencing/owner/IS DISTINCT FROM guard (RETURNING fact_id yields 0 rows).
	rec := &recordingExecQueryer{queryRows: []db.Rows{&stubRows{}}}
	stream := make(chan factmeta.Envelope, 1)
	stream <- factmeta.Envelope{
		FactID:       "suppression_fact_filtered",
		ScopeID:      vulnerabilitySuppressionScopeID,
		GenerationID: "suppression_gen_1",
		FactKind:     factmeta.VulnerabilitySuppressionFactKind,
		ObservedAt:   time.Date(2026, 4, 15, 15, 0, 0, 0, time.UTC),
		SourceRef:    factmeta.Ref{SourceSystem: "eshu_policy", FactKey: "supp-1"},
	}
	close(stream)

	stats, err := upsertStreamingFacts(
		context.Background(), rec, stream,
		vulnerabilitySuppressionScopeID, "suppression_gen_1", nil,
	)
	if err != nil {
		t.Fatalf("upsertStreamingFacts error: %v", err)
	}
	if stats.Rows != 0 || stats.Batches != 0 {
		t.Fatalf("stats = %+v, want {Rows:0 Batches:0}", stats)
	}
}

func TestProjectorQueueEnqueueParityAndNotify(t *testing.T) {
	t.Parallel()

	loc := time.FixedZone("EST", -5*3600)
	nowLocal := time.Date(2026, 4, 15, 11, 0, 0, 0, loc)
	wantUTC := nowLocal.UTC()

	t.Run("inserted row emits projector wake notify", func(t *testing.T) {
		t.Parallel()
		rec := &recordingExecQueryer{
			execResults: []sql.Result{
				stubSQLResult{rowsAffected: 1},
				stubSQLResult{rowsAffected: 1},
			},
		}
		q := ProjectorQueue{database: rec, Now: func() time.Time { return nowLocal }}
		if err := q.Enqueue(context.Background(), vulnerabilitySuppressionScopeID, "suppression_gen_1"); err != nil {
			t.Fatalf("Enqueue error: %v", err)
		}
		if len(rec.calls) != 2 {
			t.Fatalf("got %d exec calls, want 2 (insert + pg_notify)", len(rec.calls))
		}

		insert := rec.calls[0]
		for _, wantCol := range []string{
			"INSERT INTO fact_work_items",
			"work_item_id", "scope_id", "generation_id", "stage", "domain", "status",
			"attempt_count", "lease_owner", "claim_until", "visible_at",
			"last_attempt_at", "next_attempt_at", "failure_class", "failure_message",
			"failure_details", "payload", "created_at", "updated_at",
			"'projector'", "'pending'", "'{}'::jsonb",
			"ON CONFLICT (work_item_id) DO NOTHING",
		} {
			if !strings.Contains(insert.query, wantCol) {
				t.Errorf("enqueueProjectorWorkQuery missing %q", wantCol)
			}
		}
		if len(insert.args) != 5 {
			t.Fatalf("insert args = %d, want 5", len(insert.args))
		}
		wantWorkItemID := "projector_" + vulnerabilitySuppressionScopeID + "_suppression_gen_1"
		if insert.args[0] != wantWorkItemID || insert.args[1] != vulnerabilitySuppressionScopeID ||
			insert.args[2] != "suppression_gen_1" || insert.args[3] != "source_local" {
			t.Errorf("insert args[0..3] = %v, want [%s %s suppression_gen_1 source_local]", insert.args[:4], wantWorkItemID, vulnerabilitySuppressionScopeID)
		}
		gotNow, ok := insert.args[4].(time.Time)
		if !ok || !gotNow.Equal(wantUTC) || gotNow.Location() != time.UTC {
			t.Errorf("insert args[4] = %v, want %v UTC", insert.args[4], wantUTC)
		}

		notify := rec.calls[1]
		if !strings.Contains(notify.query, "pg_notify($1, '')") {
			t.Errorf("notify SQL = %q, want pg_notify($1, '')", notify.query)
		}
		if len(notify.args) != 1 || notify.args[0] != wake.ChannelProjector {
			t.Errorf("notify args = %v, want [%s]", notify.args, wake.ChannelProjector)
		}
	})

	t.Run("conflict no-op skips projector wake notify", func(t *testing.T) {
		t.Parallel()
		rec := &recordingExecQueryer{
			execResults: []sql.Result{stubSQLResult{rowsAffected: 0}},
		}
		q := ProjectorQueue{database: rec, Now: func() time.Time { return nowLocal }}
		if err := q.Enqueue(context.Background(), vulnerabilitySuppressionScopeID, "suppression_gen_1"); err != nil {
			t.Fatalf("Enqueue error: %v", err)
		}
		if len(rec.calls) != 1 {
			t.Fatalf("got %d exec calls on conflict, want 1 (no pg_notify)", len(rec.calls))
		}
	})

	t.Run("validation and error propagation", func(t *testing.T) {
		t.Parallel()
		if err := (ProjectorQueue{}).Enqueue(context.Background(), "s", "g"); err == nil {
			t.Error("nil database: expected error")
		}
		if err := (ProjectorQueue{database: &recordingExecQueryer{}}).Enqueue(context.Background(), "", "g"); err == nil {
			t.Error("empty scopeID: expected error")
		}
		if err := (ProjectorQueue{database: &recordingExecQueryer{}}).Enqueue(context.Background(), "s", ""); err == nil {
			t.Error("empty generationID: expected error")
		}
		notifyErr := errors.New("notify boom")
		rec := &recordingExecQueryer{
			execResults: []sql.Result{stubSQLResult{rowsAffected: 1}},
			execErrs:    []error{nil, notifyErr},
		}
		q := ProjectorQueue{database: rec}
		if err := q.Enqueue(context.Background(), "s", "g"); !errors.Is(err, notifyErr) {
			t.Errorf("notify error = %v, want wrapping %v", err, notifyErr)
		}
	})
}

func TestReducerQueueEnqueueBatchCTEParity(t *testing.T) {
	t.Parallel()

	rec := &recordingExecQueryer{
		execResults: []sql.Result{stubSQLResult{rowsAffected: 1}},
	}
	now := time.Date(2026, 4, 15, 16, 0, 0, 0, time.UTC)
	q := NewReducerQueue(rec, "owner-1", time.Minute)
	inserted, err := q.enqueueReducerBatch(context.Background(), []ReducerIntent{{
		ScopeID:      "holder-scope-1",
		GenerationID: "gen-1",
		Domain:       DomainSupplyChainImpact,
		EntityKey:    "supply_chain_impact:holder-scope-1",
		Reason:       "re-derive",
		SourceSystem: "reducer",
		Payload:      map[string]any{"k": "v"},
	}}, now)
	if err != nil {
		t.Fatalf("enqueueReducerBatch error: %v", err)
	}
	if inserted != 1 {
		t.Fatalf("inserted = %d, want 1", inserted)
	}
	if len(rec.calls) != 1 {
		t.Fatalf("got %d exec calls, want 1", len(rec.calls))
	}
	sqlText := rec.calls[0].query
	wantFence := "SELECT pg_advisory_xact_lock_shared(hashtext('" + lockstore.ReducerWorkItemScopeFenceLockNamespace + "'), hashtext(ordered_scopes.scope_id))"
	for _, want := range []string{
		"WITH ordered_scopes AS MATERIALIZED",
		wantFence,
		"FROM ordered_scopes",
		"INSERT INTO fact_work_items",
		"ON CONFLICT (work_item_id) DO NOTHING",
	} {
		if !strings.Contains(sqlText, want) {
			t.Errorf("enqueueReducerBatch SQL missing %q;\ngot:\n%s", want, sqlText)
		}
	}
}
