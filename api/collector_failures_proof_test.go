// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/eshu-hq/eshu-api/internal/adminread"
)

// errFailuresProofShape fails a Scan the proof pool did not stage for.
var errFailuresProofShape = errors.New("collector-failures proof pool: scan shape mismatch")

// failuresProofRows serves staged records behind pgx.Rows for the
// production adminread reader; nil scans as SQL NULL.
type failuresProofRows struct {
	records [][]any
	pos     int
}

func (r *failuresProofRows) Next() bool { return r.pos < len(r.records) }

func (r *failuresProofRows) Scan(dest ...any) error {
	if r.pos >= len(r.records) || len(dest) != len(r.records[r.pos]) {
		return errFailuresProofShape
	}
	rec := r.records[r.pos]
	r.pos++
	for i, value := range rec {
		target := reflect.ValueOf(dest[i]).Elem()
		switch {
		case value == nil:
			target.SetZero()
		case reflect.TypeOf(value).AssignableTo(target.Type()):
			target.Set(reflect.ValueOf(value))
		case target.Kind() == reflect.Pointer:
			ptr := reflect.New(target.Type().Elem())
			ptr.Elem().Set(reflect.ValueOf(value))
			target.Set(ptr)
		default:
			return errFailuresProofShape
		}
	}
	return nil
}

func (r *failuresProofRows) Err() error                                   { return nil }
func (r *failuresProofRows) Close()                                       {}
func (r *failuresProofRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *failuresProofRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *failuresProofRows) Values() ([]any, error)                       { return nil, nil }
func (r *failuresProofRows) RawValues() [][]byte                          { return nil }
func (r *failuresProofRows) Conn() *pgx.Conn                              { return nil }
func (r *failuresProofRows) TypeMap() *pgtype.Map                         { return nil }

// failuresProofPool answers the three statements by shape: a primary,
// one projected enabled instance, and one failure. It emits no spans
// by design.
type failuresProofPool struct{}

func (failuresProofPool) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	switch {
	case strings.Contains(sql, "pg_is_in_recovery"):
		return &failuresProofRows{records: [][]any{{false}}}, nil
	case strings.Contains(sql, "FROM collector_instances"):
		return &failuresProofRows{records: [][]any{{true, nil, false, nil, true}}}, nil
	default:
		at := time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC)
		return &failuresProofRows{records: [][]any{{"s1", "permission_hidden", "fetch_page", at, "w1", false, nil}}}, nil
	}
}

func (failuresProofPool) Close() {}

// TestCollectorFailuresProofRead is the P-READ proof: the shared-key ON
// success emits the reader's three postgresql/read spans from the
// production store path (the pool emits none), the credential-less
// denial stays span-silent, and every leg has zero core-origin calls.
func TestCollectorFailuresProofRead(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey).WithCollectorFailuresCompute(true).
		WithCollectorFailureStore(adminread.NewStoreFromPool(failuresProofPool{}))
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "collector-failures local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: adminCollectorFailuresQueryPath, Credential: "valid", Body: collectorFailuresBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 3, Max: 3}},
		},
		{
			Name: "collector-failures denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: adminCollectorFailuresQueryPath, Credential: "missing", Body: collectorFailuresBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestCollectorFailuresProofFlow is the P-FLOW proof: an ordered
// shared-key flow (field 400, success, v1-alias success) with zero core
// calls and the six store spans of the two reads, plus the denial case.
func TestCollectorFailuresProofFlow(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey).WithCollectorFailuresCompute(true).
		WithCollectorFailureStore(adminread.NewStoreFromPool(failuresProofPool{}))
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "collector-failures ordered flow", Kind: ProofFlow,
			Requests: []ProofRequest{
				{Method: http.MethodPost, Path: adminCollectorFailuresQueryPath, Credential: "valid", Body: `{}`},
				{Method: http.MethodPost, Path: adminCollectorFailuresQueryPath, Credential: "valid", Body: collectorFailuresBody},
				{Method: http.MethodPost, Path: "/api/v1/admin/collector-failures/query", Credential: "valid", Body: collectorFailuresBody},
			},
			WantStatuses: []int{http.StatusBadRequest, http.StatusOK, http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 6, Max: 6}},
		},
		{
			Name: "collector-failures flow denial", Kind: ProofFlow,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: adminCollectorFailuresQueryPath + "/", Credential: "missing", Body: collectorFailuresBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
