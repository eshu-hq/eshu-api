// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"unsafe"

	"github.com/jackc/pgx/v5/pgconn"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// deltaUnionUpstreamFile is the byte-exact core copy at the
// go/apilib/v0.4.0 tag commit (725b5a89), gated by
// scripts/check-parity.sh.
const deltaUnionUpstreamFile = "../../contracts/upstream/delta_union_completeness_postgres.go"

// TestDeltaUnionSQLMatchesUpstream parses the pinned core reader and
// proves the four statements here are byte-identical to the core
// constants: the satellite reproduces the core reads, it never
// rewrites them.
func TestDeltaUnionSQLMatchesUpstream(t *testing.T) {
	t.Parallel()

	file, err := parser.ParseFile(token.NewFileSet(), filepath.Clean(deltaUnionUpstreamFile), nil, 0)
	if err != nil {
		t.Fatalf("parse upstream copy: %v", err)
	}
	upstream := map[string]string{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok {
					continue
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatalf("unquote %s: %v", name.Name, err)
				}
				upstream[name.Name] = value
			}
		}
	}
	for name, local := range map[string]string{
		"deltaUnionActiveGenerationsQuery": deltaUnionActiveGenerationsQuery,
		"deltaUnionActiveBaseQuery":        deltaUnionActiveBaseQuery,
		"deltaUnionActiveFactsQuery":       deltaUnionActiveFactsQuery,
		"deltaUnionActiveDeltaRepoQuery":   deltaUnionActiveDeltaRepoQuery,
	} {
		want, ok := upstream[name]
		if !ok {
			t.Errorf("upstream copy has no constant %s", name)
			continue
		}
		if local != want {
			t.Errorf("%s drifted from the core constant:\n got %q\nwant %q", name, local, want)
		}
	}
}

// TestDeltaUnionReadFlowParity drives the core flow over a fake pool:
// primary check, active generations, base resolution for the delta,
// facts for both generations, then the delta's repository paths. Rows
// without a repo_id drop, repo_id is trimmed, and malformed path JSON
// is ignored exactly as core ignores it.
func TestDeltaUnionReadFlowParity(t *testing.T) {
	t.Parallel()

	pool := &deltaFakePool{
		actives: [][]any{
			{"s1", "g-delta", true, " c-base "},
			{"s2", "g-full", false, ""},
		},
		bases: [][]any{{"s1", "g-base"}},
		facts: [][]any{
			factRecord("s1", " repo-1 ", "g-delta", "active", true, "file", "k1", "a.go", false, false),
			factRecord("s1", nil, "g-delta", "active", true, "file", "k2", "b.go", false, false),
			factRecord("s1", "  ", "g-delta", "active", true, "file", "k3", "c.go", false, false),
			factRecord("s1", "repo-1", "g-base", "superseded", false, "content_entity", "k4", "a.go", false, true),
			factRecord("s2", "repo-2", "g-full", "active", false, "file", "k5", "z.go", true, false),
		},
		deltas: [][]any{{"s1", `["a.go"]`, `not-json`}},
	}
	store := NewStoreFromPool(pool)
	ctx, rec := withDeltaRecorder(context.Background())

	snap, err := store.ReadDeltaUnionActive(ctx, []string{"s1", "s2"})
	if err != nil {
		t.Fatalf("ReadDeltaUnionActive: %v", err)
	}
	wantStatements := []string{
		deltaUnionPrimaryQuery,
		deltaUnionActiveGenerationsQuery,
		deltaUnionActiveBaseQuery,
		deltaUnionActiveFactsQuery,
		deltaUnionActiveDeltaRepoQuery,
	}
	if got := pool.statements(); !reflect.DeepEqual(got, wantStatements) {
		t.Fatalf("statements = %q, want %q", got, wantStatements)
	}
	// Argument parity with core: ($1 = len==0, $2 = filter), then the
	// trimmed baseline, then the wanted pairs in actives-then-bases
	// order, then the delta scopes and their active generations.
	if got := pool.calls[1].args; !reflect.DeepEqual(got, []any{false, []string{"s1", "s2"}}) {
		t.Errorf("active args = %#v", got)
	}
	if got := pool.calls[2].args; !reflect.DeepEqual(got, []any{[]string{"s1"}, []string{"c-base"}}) {
		t.Errorf("base args = %#v", got)
	}
	if got := pool.calls[3].args; !reflect.DeepEqual(got, []any{[]string{"s1", "s2", "s1"}, []string{"g-delta", "g-full", "g-base"}}) {
		t.Errorf("facts args = %#v", got)
	}
	if got := pool.calls[4].args; !reflect.DeepEqual(got, []any{[]string{"s1"}, []string{"g-delta"}}) {
		t.Errorf("delta args = %#v", got)
	}
	wantRows := []apilibadmin.DeltaUnionActiveRow{
		{RepoID: "repo-1", ScopeID: "s1", GenerationID: "g-delta", GenerationStatus: "active", IsDelta: true, Kind: "file", StableKey: "k1", Path: "a.go"},
		{RepoID: "repo-1", ScopeID: "s1", GenerationID: "g-base", GenerationStatus: "superseded", Kind: "content_entity", StableKey: "k4", Path: "a.go", Entity: true},
		{RepoID: "repo-2", ScopeID: "s2", GenerationID: "g-full", GenerationStatus: "active", Kind: "file", StableKey: "k5", Path: "z.go", Tombstone: true},
	}
	if !reflect.DeepEqual(snap.Rows, wantRows) {
		t.Errorf("rows = %#v\nwant %#v", snap.Rows, wantRows)
	}
	wantDeltas := map[string]apilibadmin.DeltaUnionDeltaPaths{
		"s1": {BaselineCommit: "c-base", Changed: []string{"a.go"}},
	}
	if !reflect.DeepEqual(snap.Deltas, wantDeltas) {
		t.Errorf("deltas = %#v, want %#v", snap.Deltas, wantDeltas)
	}
	spans := rec.Snapshot()
	if len(spans) != 5 {
		t.Fatalf("spans = %d, want one per statement (5): %v", len(spans), spans)
	}
	for _, span := range spans {
		if span.System != storespans.StoreSystemPostgreSQL || span.Operation != storespans.StoreOpRead {
			t.Errorf("span %+v is not a postgresql read", span)
		}
	}
}

// TestDeltaUnionReadInternsStrings pins the memory guard: repeated
// scope, repo, generation, status, kind, and path values share one
// backing string across rows.
func TestDeltaUnionReadInternsStrings(t *testing.T) {
	t.Parallel()

	pool := &deltaFakePool{
		actives: [][]any{{"s1", "g1", false, ""}},
		facts: [][]any{
			factRecord("s1", "r1", "g1", "active", false, "file", "k1", "a.go", false, false),
			factRecord("s1", "r1", "g1", "active", false, "file", "k2", "a.go", false, false),
		},
	}
	snap, err := NewStoreFromPool(pool).ReadDeltaUnionActive(context.Background(), []string{"s1"})
	if err != nil {
		t.Fatalf("ReadDeltaUnionActive: %v", err)
	}
	if len(snap.Rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(snap.Rows))
	}
	a, b := snap.Rows[0], snap.Rows[1]
	for name, pair := range map[string][2]string{
		"scope": {a.ScopeID, b.ScopeID}, "repo": {a.RepoID, b.RepoID},
		"generation": {a.GenerationID, b.GenerationID}, "status": {a.GenerationStatus, b.GenerationStatus},
		"kind": {a.Kind, b.Kind}, "path": {a.Path, b.Path},
	} {
		if unsafe.StringData(pair[0]) != unsafe.StringData(pair[1]) {
			t.Errorf("%s strings are not interned", name)
		}
	}
}

// TestDeltaUnionReadNoActives answers an empty snapshot after the
// primary check and the active read: no facts query runs.
func TestDeltaUnionReadNoActives(t *testing.T) {
	t.Parallel()

	pool := &deltaFakePool{}
	snap, err := NewStoreFromPool(pool).ReadDeltaUnionActive(context.Background(), []string{"unknown"})
	if err != nil {
		t.Fatalf("ReadDeltaUnionActive: %v", err)
	}
	if len(snap.Rows) != 0 || len(snap.Deltas) != 0 || snap.Deltas == nil {
		t.Errorf("snapshot = %#v, want empty rows and an empty non-nil delta map", snap)
	}
	if got := len(pool.statements()); got != 2 {
		t.Errorf("statements = %d, want 2 (primary + actives)", got)
	}
}

// TestDeltaUnionReadRefusesEmptyFilter pins the fleet guard: an empty
// or all-blank filter never reaches the database, so the core
// `$1 = true` fleet read can never run here.
func TestDeltaUnionReadRefusesEmptyFilter(t *testing.T) {
	t.Parallel()

	for _, filter := range [][]string{nil, {}, {"", "  "}} {
		pool := &deltaFakePool{}
		_, err := NewStoreFromPool(pool).ReadDeltaUnionActive(context.Background(), filter)
		if !errors.Is(err, apilibadmin.ErrDeltaUnionScopeRequired) {
			t.Errorf("filter %q: err = %v, want ErrDeltaUnionScopeRequired", filter, err)
		}
		if n := len(pool.statements()); n != 0 {
			t.Errorf("filter %q: statements = %d, want 0", filter, n)
		}
	}
}

// TestDeltaUnionReadRefusesReplica pins the primary-only contract: a
// hot standby answers the typed unconfigured error after the single
// recovery probe.
func TestDeltaUnionReadRefusesReplica(t *testing.T) {
	t.Parallel()

	pool := &deltaFakePool{inRecov: true}
	_, err := NewStoreFromPool(pool).ReadDeltaUnionActive(context.Background(), []string{"s1"})
	if !errors.Is(err, ErrDeltaUnionReplica) {
		t.Fatalf("err = %v, want ErrDeltaUnionReplica", err)
	}
	var unconfigured interface{ DeltaUnionUnconfigured() bool }
	if !errors.As(err, &unconfigured) || !unconfigured.DeltaUnionUnconfigured() {
		t.Errorf("err = %v does not report DeltaUnionUnconfigured", err)
	}
	assertDeltaStep(t, err, DeltaUnionStepPrimary, "")
	if got := pool.statements(); !reflect.DeepEqual(got, []string{deltaUnionPrimaryQuery}) {
		t.Errorf("statements = %q, want only the recovery probe", got)
	}
}

// TestDeltaUnionReadMapsTheNotPrimaryPinToReplica pins the connect-time
// pin mapping: a standby refusal from the pooler (adminwrite.ErrNotPrimary
// on the primary probe) is the same verdict as an in-recovery answer —
// the permanent unconfigured 503 at the primary step.
func TestDeltaUnionReadMapsTheNotPrimaryPinToReplica(t *testing.T) {
	t.Parallel()

	pool := &deltaFakePool{queryErr: map[string]error{
		deltaUnionPrimaryQuery: fmt.Errorf("connect: %w", adminwrite.ErrNotPrimary),
	}}
	_, err := NewStoreFromPool(pool).ReadDeltaUnionActive(context.Background(), []string{"s1"})
	if !errors.Is(err, ErrDeltaUnionReplica) {
		t.Fatalf("err = %v, want ErrDeltaUnionReplica", err)
	}
	var unconfigured interface{ DeltaUnionUnconfigured() bool }
	if !errors.As(err, &unconfigured) || !unconfigured.DeltaUnionUnconfigured() {
		t.Errorf("err = %v does not report DeltaUnionUnconfigured", err)
	}
	assertDeltaStep(t, err, DeltaUnionStepPrimary, "")
	if got := pool.statements(); !reflect.DeepEqual(got, []string{deltaUnionPrimaryQuery}) {
		t.Errorf("statements = %q, want only the recovery probe", got)
	}
}

// TestDeltaUnionReadFactRowCap pins the memory bound: one row past the
// cap aborts the scan with the narrow-the-filter cap error, and no
// delta-path read runs after it.
func TestDeltaUnionReadFactRowCap(t *testing.T) {
	t.Parallel()

	pool := &deltaFakePool{
		actives: [][]any{{"s1", "g1", false, ""}},
		facts: [][]any{
			factRecord("s1", "r", "g1", "active", false, "file", "k1", "a", false, false),
			factRecord("s1", "r", "g1", "active", false, "file", "k2", "b", false, false),
			factRecord("s1", "r", "g1", "active", false, "file", "k3", "c", false, false),
		},
	}
	store := NewStoreFromPool(pool)
	store.deltaUnionFactRowCap = 2
	_, err := store.ReadDeltaUnionActive(context.Background(), []string{"s1"})
	var capErr *apilibadmin.DeltaUnionCapError
	if !errors.As(err, &capErr) {
		t.Fatalf("err = %v, want *DeltaUnionCapError", err)
	}
	if capErr.Count != 3 || capErr.Limit != 2 || capErr.Unit != DeltaUnionFactRowCapUnit {
		t.Errorf("cap error = %+v, want {3 2 %q}", capErr, DeltaUnionFactRowCapUnit)
	}
	want := "delta union completeness covers 3 or more fact rows, past the 2 cap: narrow the scope filter"
	if capErr.Error() != want {
		t.Errorf("cap text = %q, want %q", capErr.Error(), want)
	}
	assertDeltaStep(t, err, DeltaUnionStepFacts, "")
}

// TestDeltaUnionReadDefaultCap pins the census-recorded default.
func TestDeltaUnionReadDefaultCap(t *testing.T) {
	t.Parallel()

	if DefaultDeltaUnionFactRowCap != 300000 {
		t.Errorf("DefaultDeltaUnionFactRowCap = %d, want 300000", DefaultDeltaUnionFactRowCap)
	}
	if got := (&Store{}).factRowCap(); got != DefaultDeltaUnionFactRowCap {
		t.Errorf("default fact-row cap = %d, want %d", got, DefaultDeltaUnionFactRowCap)
	}
}

// TestDeltaUnionReadErrorsCarryStepAndSQLState pins the typed error for
// every statement: query and iteration failures carry the closed step
// label, the SQLSTATE when the server sent one, and unwrap to the
// cause.
func TestDeltaUnionReadErrorsCarryStepAndSQLState(t *testing.T) {
	t.Parallel()

	pgErr := &pgconn.PgError{Code: "42501", Message: "permission denied for table fact_records secret-detail"}
	base := func() *deltaFakePool {
		return &deltaFakePool{
			actives: [][]any{{"s1", "g1", true, "c1"}},
			bases:   [][]any{{"s1", "g0"}},
			facts:   [][]any{factRecord("s1", "r", "g1", "active", true, "file", "k", "a", false, false)},
			deltas:  [][]any{{"s1", `[]`, `[]`}},
		}
	}
	for _, tc := range []struct {
		statement string
		step      string
		viaRows   bool
	}{
		{deltaUnionPrimaryQuery, DeltaUnionStepPrimary, false},
		{deltaUnionActiveGenerationsQuery, DeltaUnionStepActiveGenerations, false},
		{deltaUnionActiveGenerationsQuery, DeltaUnionStepActiveGenerations, true},
		{deltaUnionActiveBaseQuery, DeltaUnionStepBaseGenerations, false},
		{deltaUnionActiveBaseQuery, DeltaUnionStepBaseGenerations, true},
		{deltaUnionActiveFactsQuery, DeltaUnionStepFacts, false},
		{deltaUnionActiveFactsQuery, DeltaUnionStepFacts, true},
		{deltaUnionActiveDeltaRepoQuery, DeltaUnionStepDeltaPaths, false},
		{deltaUnionActiveDeltaRepoQuery, DeltaUnionStepDeltaPaths, true},
	} {
		pool := base()
		if tc.viaRows {
			pool.rowsErr = map[string]error{tc.statement: pgErr}
		} else {
			pool.queryErr = map[string]error{tc.statement: pgErr}
		}
		_, err := NewStoreFromPool(pool).ReadDeltaUnionActive(context.Background(), []string{"s1"})
		if !errors.Is(err, pgErr) {
			t.Errorf("%s rows=%v: err = %v, want it to wrap the pg error", tc.step, tc.viaRows, err)
			continue
		}
		assertDeltaStep(t, err, tc.step, "42501")
	}
}

// TestDeltaUnionReadScanShapeFailure pins that a scan failure on every
// statement surfaces as the typed step error.
func TestDeltaUnionReadScanShapeFailure(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		pool *deltaFakePool
		step string
	}{
		{"primary", &deltaFakePool{primary: [][]any{{"not-a-bool"}}}, DeltaUnionStepPrimary},
		{"actives", &deltaFakePool{actives: [][]any{{"s1"}}}, DeltaUnionStepActiveGenerations},
		{"bases", &deltaFakePool{actives: [][]any{{"s1", "g1", true, "c"}}, bases: [][]any{{"s1"}}}, DeltaUnionStepBaseGenerations},
		{"facts", &deltaFakePool{actives: [][]any{{"s1", "g1", false, ""}}, facts: [][]any{{"s1"}}}, DeltaUnionStepFacts},
		{"deltas", &deltaFakePool{actives: [][]any{{"s1", "g1", true, "c"}}, deltas: [][]any{{"s1"}}}, DeltaUnionStepDeltaPaths},
	} {
		store := NewStoreFromPool(tc.pool)
		_, err := store.ReadDeltaUnionActive(context.Background(), []string{"s1"})
		if !errors.Is(err, errDeltaFakeShape) {
			t.Errorf("%s: err = %v, want the scan failure", tc.name, err)
			continue
		}
		assertDeltaStep(t, err, tc.step, "")
	}
}

// TestDeltaUnionReadPreservesContextErrors pins that cancel and
// deadline failures stay visible through the typed error, so the route
// answers 499 for a caller cancel and the fixed 500 for a deadline.
func TestDeltaUnionReadPreservesContextErrors(t *testing.T) {
	t.Parallel()

	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		pool := &deltaFakePool{
			actives:  [][]any{{"s1", "g1", false, ""}},
			queryErr: map[string]error{deltaUnionActiveFactsQuery: cause},
		}
		_, err := NewStoreFromPool(pool).ReadDeltaUnionActive(context.Background(), []string{"s1"})
		if !errors.Is(err, cause) {
			t.Errorf("cause %v: err = %v does not unwrap to it", cause, err)
		}
		assertDeltaStep(t, err, DeltaUnionStepFacts, "")
	}
}

// TestDeltaUnionReadNilStore fails closed without a pool.
func TestDeltaUnionReadNilStore(t *testing.T) {
	t.Parallel()

	var nilStore *Store
	if _, err := nilStore.ReadDeltaUnionActive(context.Background(), []string{"s1"}); err == nil {
		t.Error("nil store: want an error")
	}
	if _, err := (&Store{}).ReadDeltaUnionActive(context.Background(), []string{"s1"}); err == nil {
		t.Error("nil pool: want an error")
	}
}

// TestDeltaUnionReadErrorText keeps the typed error text free of
// anything but the step, the SQLSTATE, and the wrapped cause.
func TestDeltaUnionReadErrorText(t *testing.T) {
	t.Parallel()

	err := &DeltaUnionReadError{Step: DeltaUnionStepFacts, SQLStateCode: "57014", Err: context.DeadlineExceeded}
	want := "adminread: read delta union facts (sqlstate 57014): context deadline exceeded"
	if err.Error() != want {
		t.Errorf("Error() = %q, want %q", err.Error(), want)
	}
	err = &DeltaUnionReadError{Step: DeltaUnionStepFacts, Err: context.Canceled}
	if err.Error() != "adminread: read delta union facts: context canceled" {
		t.Errorf("Error() = %q", err.Error())
	}
	if err.DeltaUnionStep() != DeltaUnionStepFacts || err.SQLState() != "" {
		t.Errorf("accessors = (%q, %q)", err.DeltaUnionStep(), err.SQLState())
	}
	if ErrDeltaUnionReplica.Error() == "" {
		t.Error("replica error text is empty")
	}
}

// assertDeltaStep checks the typed step label and SQLSTATE on err.
func assertDeltaStep(t *testing.T, err error, step, sqlstate string) {
	t.Helper()
	var typed *DeltaUnionReadError
	if !errors.As(err, &typed) {
		t.Fatalf("err = %v, want *DeltaUnionReadError", err)
	}
	if typed.DeltaUnionStep() != step || typed.SQLState() != sqlstate {
		t.Errorf("step/sqlstate = (%q, %q), want (%q, %q)", typed.DeltaUnionStep(), typed.SQLState(), step, sqlstate)
	}
}

// withDeltaRecorder attaches an in-memory span recorder to ctx.
func withDeltaRecorder(ctx context.Context) (context.Context, *storespans.RecordingStoreSpans) {
	rec := &storespans.RecordingStoreSpans{}
	return storespans.WithStoreSpanRecorder(ctx, rec), rec
}
