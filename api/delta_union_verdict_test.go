// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// deltaUnionUpstreamHandler is the byte-exact core route copy at the
// go/apilib/v0.4.0 tag commit (725b5a89), gated by check-parity.sh.
const deltaUnionUpstreamHandler = "../contracts/upstream/delta_union_completeness_handler.go"

// fakeReplicaErr mimics the adminread primary-only refusal by method.
type fakeReplicaErr struct{}

func (fakeReplicaErr) Error() string                { return "replica hunter2" }
func (fakeReplicaErr) DeltaUnionUnconfigured() bool { return true }

// fakeStepErr mimics the adminread typed step error by method.
type fakeStepErr struct {
	step, sqlstate string
	err            error
}

func (e fakeStepErr) Error() string          { return "step " + e.step + " hunter2: " + e.err.Error() }
func (e fakeStepErr) Unwrap() error          { return e.err }
func (e fakeStepErr) DeltaUnionStep() string { return e.step }
func (e fakeStepErr) SQLState() string       { return e.sqlstate }

// fakeGraphErr mimics the graphread typed error by method.
type fakeGraphErr struct {
	sentinel     error
	reason, code string
}

func (e fakeGraphErr) Error() string           { return "graph hunter2" }
func (e fakeGraphErr) Unwrap() error           { return e.sentinel }
func (e fakeGraphErr) GraphReason() string     { return e.reason }
func (e fakeGraphErr) GraphStatusCode() string { return e.code }

// TestDeltaUnionVerdictMatrix pins every store-failure answer in both
// negotiated shapes: core {status,detail} for the non-verdict classes
// regardless of Accept, the apilib graph verdicts (plain and envelope),
// Retry-After only on the retryable 503, and no backend text anywhere.
func TestDeltaUnionVerdictMatrix(t *testing.T) {
	t.Parallel()

	rowCap := fakeStepErr{step: "facts", err: &apilibadmin.DeltaUnionCapError{Count: 300001, Limit: 300000, Unit: "fact rows", AtLeast: true}}
	for _, tc := range []struct {
		name       string
		err        error
		status     int
		plain      string
		envelope   string
		retryAfter bool
	}{
		{
			"row cap", fmt.Errorf("read delta union active: %w", rowCap), http.StatusInternalServerError,
			`{"detail":"delta union completeness covers at least 300001 fact rows, past the 300000 cap: narrow the scope filter","status":"error"}` + "\n", "", false,
		},
		{
			"repo cap", &apilibadmin.DeltaUnionCapError{Count: 501, Limit: 500, Unit: "repositories"}, http.StatusInternalServerError,
			`{"detail":"delta union completeness covers 501 repositories, past the 500 cap: narrow the scope filter","status":"error"}` + "\n", "", false,
		},
		{
			"pg failure",
			fakeStepErr{step: "facts", sqlstate: "42501", err: errors.New("permission denied")},
			http.StatusInternalServerError,
			`{"detail":"delta-union completeness check failed","status":"error"}` + "\n", "", false,
		},
		{
			"pg deadline",
			fakeStepErr{step: "facts", sqlstate: "57014", err: context.DeadlineExceeded},
			http.StatusInternalServerError,
			`{"detail":"delta-union completeness check failed","status":"error"}` + "\n", "", false,
		},
		{
			"replica", fmt.Errorf("wrapped: %w", fakeReplicaErr{}), http.StatusServiceUnavailable,
			`{"detail":"The delta-union completeness check is not configured on this API instance.","status":"unavailable"}` + "\n", "", false,
		},
		{
			"graph unavailable",
			fakeGraphErr{sentinel: apilibadmin.ErrGraphUnavailable, reason: "connectivity"},
			http.StatusServiceUnavailable,
			`{"detail":"graph temporarily unavailable; retry after graph health is restored","status":"error"}` + "\n",
			`{"data":null,"truth":null,"error":{"code":"backend_unavailable","message":"graph temporarily unavailable; retry after graph health is restored","capability":"operator.delta_union_completeness.check"}}` + "\n", true,
		},
		{
			"graph deadline",
			fakeGraphErr{sentinel: apilibadmin.ErrGraphReadDeadline, reason: "deadline", code: "Neo.ClientError.Transaction.TransactionTimedOut"},
			http.StatusGatewayTimeout,
			`{"detail":"graph query exceeded its deadline","status":"error"}` + "\n",
			`{"data":null,"truth":null,"error":{"code":"backend_timeout","message":"graph query exceeded its deadline","capability":"operator.delta_union_completeness.check"}}` + "\n", false,
		},
		{
			"snapshot refused", apilibadmin.ErrSnapshotExportRefused, http.StatusServiceUnavailable,
			`{"detail":"shared-snapshot read refused: the PostgreSQL reader build is not qualified for snapshot export","status":"error"}` + "\n",
			`{"data":null,"truth":null,"error":{"code":"backend_unavailable","message":"shared-snapshot read refused: the PostgreSQL reader build is not qualified for snapshot export","capability":"operator.delta_union_completeness.check","details":{"reason":"snapshot_export_unqualified"}}}` + "\n", false,
		},
		{
			"inner cancel on a live request", fmt.Errorf("x: %w", context.Canceled), http.StatusInternalServerError,
			`{"detail":"delta-union completeness check failed","status":"error"}` + "\n", "", false,
		},
	} {
		for _, accept := range []string{"application/json", EnvelopeMIME} {
			store := &fakeDeltaUnionStore{err: tc.err}
			_, handler, core := deltaUnionServer(t, store, nil)
			rec := serveDeltaUnion(handler, "/api/v0/admin/delta-union/completeness?scope=s1", accept)
			want := tc.plain
			if accept == EnvelopeMIME && tc.envelope != "" {
				want = tc.envelope
			}
			if rec.Code != tc.status || rec.Body.String() != want {
				t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.name, accept, rec.Code, rec.Body.String(), tc.status, want)
			}
			if got := rec.Header().Get("Retry-After") != ""; got != tc.retryAfter {
				t.Errorf("%s Accept %q: Retry-After present = %v, want %v", tc.name, accept, got, tc.retryAfter)
			}
			if tc.retryAfter && rec.Header().Get("Retry-After") != "2" {
				t.Errorf("%s: Retry-After = %q, want 2", tc.name, rec.Header().Get("Retry-After"))
			}
			if strings.Contains(rec.Body.String(), "hunter2") || core.hits != 0 {
				t.Errorf("%s: backend text leaked or core contacted (hits %d)", tc.name, core.hits)
			}
		}
	}
}

// TestDeltaUnionClientCancelAnswers499 pins the core client-cancel
// mapping: the request context is canceled and the error wraps
// context.Canceled, so the hook answers 499 with the fixed text.
func TestDeltaUnionClientCancelAnswers499(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := authedRequest(http.MethodGet, "/api/v0/admin/delta-union/completeness?scope=s1").WithContext(ctx)
	rec := httptest.NewRecorder()
	if !deltaUnionStoreError(rec, req, fakeStepErr{step: "facts", err: context.Canceled}) {
		t.Fatal("hook did not claim the error")
	}
	if rec.Code != 499 || rec.Body.String() != `{"detail":"delta-union completeness check failed","status":"error"}`+"\n" {
		t.Errorf("cancel = %d %q, want 499 with the fixed text", rec.Code, rec.Body.String())
	}
}

// TestDeltaUnionPaddedScopeDivergence pins named divergence 5a: the
// apilib handler trims each scope before the check, so the ON lane
// answers for "s1" where core passes " s1 " through and reports the
// padded scope skipped. Accepted: the trimmed answer is the accurate
// one; the census names it.
func TestDeltaUnionPaddedScopeDivergence(t *testing.T) {
	t.Parallel()

	store := &fakeDeltaUnionStore{report: deltaUnionTestReport()}
	_, handler, _ := deltaUnionServer(t, store, nil)
	rec := serveDeltaUnion(handler, "/api/v0/admin/delta-union/completeness?scope=%20s1%20&scope=s2", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if len(store.scopes) != 1 || strings.Join(store.scopes[0], ",") != "s1,s2" {
		t.Errorf("store scopes = %q, want the trimmed [s1 s2] (core would pass \" s1 \")", store.scopes)
	}
}

// TestDeltaUnionShapesMatchUpstream derives the shape strings from the
// pinned core route copy and the pinned apilib checker, so a core text
// change at a re-pin fails here instead of drifting silently.
func TestDeltaUnionShapesMatchUpstream(t *testing.T) {
	t.Parallel()

	file, err := parser.ParseFile(token.NewFileSet(), deltaUnionUpstreamHandler, nil, 0)
	if err != nil {
		t.Fatalf("parse upstream route copy: %v", err)
	}
	literals := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if v, err := strconv.Unquote(lit.Value); err == nil {
				literals[v] = true
			}
		}
		return true
	})
	for _, want := range []string{deltaUnionUnconfiguredDetail, "unavailable", "error", "status", "detail"} {
		if !literals[want] {
			t.Errorf("core route copy has no literal %q", want)
		}
	}
	_, err = (&apilibadmin.DeltaUnionCompletenessChecker{Active: nopActive{}, Graph: nopGraph{}}).Check(context.Background(), nil)
	if err == nil || err.Error() != deltaUnionScopeRequiredDetail {
		t.Errorf("checker scope-required text = %v, want %q (core answers err.Error())", err, deltaUnionScopeRequiredDetail)
	}
	// The fixed failure text is core's deltaUnionCompletenessFailedMessage
	// (go/internal/query/admin/server_failure.go:57 at 725b5a89), which
	// apilib mirrors; a direct store error through the bare apilib path
	// exposes it.
	rec := httptest.NewRecorder()
	apilibadmin.ServeDeltaUnionCompleteness(rec, httptest.NewRequest(http.MethodGet, "/x?scope=s", nil), &fakeDeltaUnionStore{err: errors.New("x")}, nil)
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["detail"] != deltaUnionFailedDetail {
		t.Errorf("apilib fixed text = %v (%v), want %q", body, err, deltaUnionFailedDetail)
	}
}

// nopActive and nopGraph satisfy the checker ports for the text probe.
type nopActive struct{}

func (nopActive) ReadDeltaUnionActive(context.Context, []string) (apilibadmin.DeltaUnionActiveSnapshot, error) {
	return apilibadmin.DeltaUnionActiveSnapshot{}, nil
}

type nopGraph struct{}

func (nopGraph) Run(context.Context, string, map[string]any) ([]map[string]any, error) {
	return nil, nil
}

// TestDeltaUnionStatusWriterDefaultsTo200 pins the sniffing shim: a
// bare Write files 200, the first WriteHeader wins, and Retry-After is
// read at header time.
func TestDeltaUnionStatusWriterDefaultsTo200(t *testing.T) {
	t.Parallel()

	sw := &deltaUnionStatusWriter{ResponseWriter: httptest.NewRecorder()}
	_, _ = sw.Write([]byte("x"))
	if sw.status != http.StatusOK || sw.retryAfter {
		t.Errorf("bare write: %d %v", sw.status, sw.retryAfter)
	}
	sw = &deltaUnionStatusWriter{ResponseWriter: httptest.NewRecorder()}
	sw.Header().Set("Retry-After", "2")
	sw.WriteHeader(http.StatusServiceUnavailable)
	sw.WriteHeader(http.StatusOK)
	if sw.status != http.StatusServiceUnavailable || !sw.retryAfter {
		t.Errorf("header: %d %v", sw.status, sw.retryAfter)
	}
}
