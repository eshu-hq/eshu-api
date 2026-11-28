// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/adminread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// errDeltaProofShape fails a Scan the proof pool did not stage for.
var errDeltaProofShape = errors.New("delta proof pool: scan shape mismatch")

// deltaProofRows serves staged records behind pgx.Rows for the
// production adminread reader.
type deltaProofRows struct {
	records [][]any
	pos     int
}

func (r *deltaProofRows) Next() bool { return r.pos < len(r.records) }

func (r *deltaProofRows) Scan(dest ...any) error {
	if r.pos >= len(r.records) || len(dest) != len(r.records[r.pos]) {
		return errDeltaProofShape
	}
	rec := r.records[r.pos]
	r.pos++
	for i, v := range rec {
		switch slot := dest[i].(type) {
		case *string:
			*slot, _ = v.(string)
		case **string:
			s, _ := v.(string)
			*slot = &s
		case *bool:
			*slot, _ = v.(bool)
		case *[]byte:
			s, _ := v.(string)
			*slot = []byte(s)
		default:
			return errDeltaProofShape
		}
	}
	return nil
}

func (r *deltaProofRows) Err() error                                   { return nil }
func (r *deltaProofRows) Close()                                       {}
func (r *deltaProofRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *deltaProofRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *deltaProofRows) Values() ([]any, error)                       { return nil, nil }
func (r *deltaProofRows) RawValues() [][]byte                          { return nil }
func (r *deltaProofRows) Conn() *pgx.Conn                              { return nil }
func (r *deltaProofRows) TypeMap() *pgtype.Map                         { return nil }

// deltaProofPool answers the five ACTIVE statements by shape: one
// delta-active scope over its base, one file fact, one repository
// fact. It emits no spans by design.
type deltaProofPool struct{}

func (deltaProofPool) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	switch {
	case strings.Contains(sql, "pg_is_in_recovery"):
		return &deltaProofRows{records: [][]any{{false}}}, nil
	case strings.Contains(sql, "WHERE status = 'active'"):
		return &deltaProofRows{records: [][]any{{"s1", "g-delta", true, "c-base"}}}, nil
	case strings.Contains(sql, "DISTINCT ON"):
		return &deltaProofRows{records: [][]any{{"s1", "g-base"}}}, nil
	case strings.Contains(sql, "delta_relative_paths"):
		return &deltaProofRows{records: [][]any{{"s1", `["a.go"]`, `[]`}}}, nil
	default:
		return &deltaProofRows{records: [][]any{
			{"s1", "repo-1", "g-delta", "active", true, "file", "file:a.go", "a.go", false, false},
		}}, nil
	}
}

func (deltaProofPool) Close() {}

// proofSession answers the allowlisted statement with the a.go file.
type proofSession struct{}

func (proofSession) Run(context.Context, string, map[string]any, time.Duration) ([]map[string]any, error) {
	return []map[string]any{{"rel": "a.go", "entities": int64(0)}}, nil
}

func (proofSession) Close(context.Context) error { return nil }

// proofSessions is a graphread.SessionFactory that never dials.
type proofSessions struct{}

func (proofSessions) NewReadSession(context.Context) graphread.Session { return proofSession{} }
func (proofSessions) Close(context.Context) error                      { return nil }

// deltaUnionProductionStore composes the real reader and the real graph
// runner through the pinned apilib checker, as cmd/eshu-api does.
func deltaUnionProductionStore(t *testing.T) apilibadmin.DeltaUnionStore {
	t.Helper()
	env := map[string]string{
		graphread.EnvURI: "bolt://graph.invalid:7687", graphread.EnvUsername: "reader",
		graphread.EnvPassword: "pw", graphread.EnvDatabase: "neo4j",
	}
	cfg, enabled, err := graphread.LoadConfig(func(k string) string { return env[k] }, graphread.RequiredBackend)
	if err != nil || !enabled {
		t.Fatalf("graph config: %v %v", enabled, err)
	}
	runner, err := graphread.NewRunner(proofSessions{}, cfg)
	if err != nil {
		t.Fatalf("runner: %v", err)
	}
	return &apilibadmin.DeltaUnionCompletenessChecker{Active: adminread.NewStoreFromPool(deltaProofPool{}), Graph: runner}
}

// TestDeltaUnionProofRead is the P-READ proof: the shared-key ON
// success emits the reader's five postgresql/read spans and the
// runner's one neo4j/read span from the production store paths (the
// fakes emit none), the credential-less denial stays span-silent, and
// every leg has zero core-origin calls.
func TestDeltaUnionProofRead(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey).WithDeltaUnionCompute(true).
		WithDeltaUnionStore(deltaUnionProductionStore(t), 2)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "delta-union local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: adminDeltaUnionPath + "?scope=s1", Credential: "valid"}},
			WantStatuses: []int{http.StatusOK},
			WantSpans: []StoreSpanExpectation{
				{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 5, Max: 5},
				{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 1, Max: 1},
			},
		},
		{
			Name: "delta-union denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: adminDeltaUnionPath + "?scope=s1", Credential: "missing"}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestDeltaUnionProofFlow is the P-FLOW proof: an ordered shared-key
// flow (validation 400, success, v1-alias success) with zero core
// calls across the whole flow and the PG spans ahead of the graph span,
// plus the denial case.
func TestDeltaUnionProofFlow(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey).WithDeltaUnionCompute(true).
		WithDeltaUnionStore(deltaUnionProductionStore(t), 2)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "delta-union ordered flow", Kind: ProofFlow,
			Requests: []ProofRequest{
				{Method: http.MethodGet, Path: adminDeltaUnionPath, Credential: "valid"},
				{Method: http.MethodGet, Path: adminDeltaUnionPath + "?scope=s1", Credential: "valid"},
				{Method: http.MethodGet, Path: "/api/v1/admin/delta-union/completeness?scope=s1", Credential: "valid"},
			},
			WantStatuses: []int{http.StatusBadRequest, http.StatusOK, http.StatusOK},
			WantSpans: []StoreSpanExpectation{
				{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 10, Max: 10},
				{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 2, Max: 2},
			},
		},
		{
			Name: "delta-union flow denial", Kind: ProofFlow,
			Requests:     []ProofRequest{{Method: http.MethodGet, Path: adminDeltaUnionPath + "/?scope=s1", Credential: "missing"}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
